//go:build unix

package disk

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const nonblockingReadFlag = syscall.O_NONBLOCK
const openLockFlag = syscall.O_NOFOLLOW

func checkLockFile(*os.File) error { return nil }

func syncDirectory(f *os.File) error { return f.Sync() }

// LockFile takes an exclusive lock that is released when the file closes.
func LockFile(f *os.File, wait bool) error {
	flags := unix.LOCK_EX
	if !wait {
		flags |= unix.LOCK_NB
	}
	return unix.Flock(int(f.Fd()), flags)
}

// UnlockFile releases a lock before the caller closes the file.
func UnlockFile(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_UN) }

// LockDir waits for an exclusive lock on the directory, shared with the
// other processes, and returns its release.
func LockDir(path string) (unlock func(), err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := LockFile(f, true); err != nil {
		f.Close()
		return nil, err
	}
	return func() { UnlockFile(f); f.Close() }, nil
}
