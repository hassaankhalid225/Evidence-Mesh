//go:build windows

package filelock

// Windows has no flock(2). The equivalent is a byte-range lock taken with LockFileEx and
// released with UnlockFileEx (Microsoft Learn, accessed 2026-12-16):
//
//   - https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-lockfileex
//     LOCKFILE_EXCLUSIVE_LOCK "requests an exclusive lock"; LOCKFILE_FAIL_IMMEDIATELY "returns
//     immediately if it is unable to acquire the requested lock. Otherwise, it waits." For a
//     handle not opened for asynchronous I/O (os.OpenFile never sets FILE_FLAG_OVERLAPPED) "this
//     call waits until the lock is granted or an error occurs, unless the
//     LOCKFILE_FAIL_IMMEDIATELY flag is specified". "Locking a region that goes beyond the
//     current end-of-file position is not an error." "If the locking process opens the file a
//     second time, it cannot access the specified region through this second handle until it
//     unlocks the region": locks belong to the handle, so two Acquire calls (two handles)
//     exclude each other even inside one process, as flock(2) does on Unix.
//   - Same page, on crashes: "If a process terminates with a portion of a file locked or closes a
//     file that has outstanding locks, the locks are unlocked by the operating system. However,
//     the time it takes for the operating system to unlock these locks depends upon available
//     system resources." So, as on Unix, a crashed holder leaves no stale lock, but the release
//     after process exit is not necessarily immediate (the cross-process test retries for that
//     reason). Release unlocks explicitly before closing, as the page recommends.
//   - https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-unlockfileex
//     "The region to unlock must correspond exactly to an existing locked region" (hence one
//     shared lockRange) and "Locks are released before the CloseHandle function is finished
//     processing."
//
// The error LockFileEx reports when LOCKFILE_FAIL_IMMEDIATELY finds the range locked is not
// named on these pages. We treat ERROR_LOCK_VIOLATION (33, "The process cannot access the file
// because another process has locked a portion of the file.",
// https://learn.microsoft.com/en-us/windows/win32/debug/system-error-codes--0-499-, accessed
// 2026-12-16) as "busy". That LockFileEx returns exactly this code is UNVERIFIED from Microsoft
// documentation; the go-windows CI job checks it (TryAcquire must report a held lock as busy, not
// as an error). Any other error is returned as an error, never as "busy".
//
// Unlike flock(2), a LockFileEx lock is mandatory for the locked bytes: other handles cannot read
// or write them. Locking the whole file would make the holder note unreadable (Holder would then
// always return ""), so the lock covers one byte far beyond the note instead. Every Acquire locks
// the same byte, so holders still exclude each other, and readers of the note are not affected.

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// Supported reports whether this platform has an exclusive file lock (here LockFileEx).
const Supported = true

// lockOffset is the start of the locked byte: 64 KiB, far beyond the holder note (Holder accepts
// at most 80 characters), so that os.ReadFile of the note never touches the locked byte.
const lockOffset = 1 << 16

// lockRange returns the OVERLAPPED structure (it carries the offset of the range, and hEvent
// must be zero for a synchronous handle) and the length of the range. Lock and unlock use the
// same range, as UnlockFileEx requires.
func lockRange() (ol *windows.Overlapped, lenLow, lenHigh uint32) {
	return &windows.Overlapped{Offset: lockOffset, OffsetHigh: 0}, 1, 0
}

func lockFile(f *os.File, wait bool) error {
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if !wait {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	ol, lo, hi := lockRange()
	err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, lo, hi, ol)
	if err != nil && !wait && errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return errBusy
	}
	return err
}

func unlockFile(f *os.File) error {
	ol, lo, hi := lockRange()
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, lo, hi, ol)
}
