package disk

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"runtime"
	"strings"

	"golang.org/x/sys/windows"
)

const nonblockingReadFlag = 0
const openLockFlag = windows.FILE_FLAG_OPEN_REPARSE_POINT

func checkLockFile(f *os.File) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return errors.New("ロックには通常のファイルを使ってください")
	}
	return nil
}

// Windows does not flush directory handles. File data is still synced before
// publishing it, but directory entry durability depends on the filesystem.
func syncDirectory(*os.File) error { return nil }

// Lock past the end of ordinary lock files. Windows enforces byte locks on
// I/O too; rules notices continue to use the file's actual data under lock.
func lockPosition() *windows.Overlapped {
	return &windows.Overlapped{OffsetHigh: 0x40000000}
}

// LockFile takes an exclusive lock that is released when the file closes.
func LockFile(f *os.File, wait bool) error {
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if !wait {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, lockPosition())
}

// UnlockFile releases a lock before the caller closes the file.
func UnlockFile(f *os.File) error {
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, lockPosition())
}

// LockDir waits for an exclusive lock on the directory, shared with the
// other processes, and returns its release. Windows cannot lock a
// directory, so a named mutex stands for it; the system releases it when
// the process ends. The name comes from the final path of the directory,
// so that every spelling of the path meets the same mutex. A mutex belongs
// to a thread, so the caller must release it on the same goroutine.
func LockDir(path string) (unlock func(), err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0)
	f.Close()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(strings.ToLower(windows.UTF16ToString(buf[:n]))))
	name, err := windows.UTF16PtrFromString(`Global\lacia-dir-` + hex.EncodeToString(sum[:16]))
	if err != nil {
		return nil, err
	}
	runtime.LockOSThread()
	mutex, err := windows.CreateMutex(nil, false, name)
	if mutex == 0 {
		runtime.UnlockOSThread()
		return nil, err
	}
	// An abandoned mutex was held by a process that ended; it is ours now.
	if event, err := windows.WaitForSingleObject(mutex, windows.INFINITE); event != windows.WAIT_OBJECT_0 && event != windows.WAIT_ABANDONED {
		windows.CloseHandle(mutex)
		runtime.UnlockOSThread()
		return nil, err
	}
	return func() {
		windows.ReleaseMutex(mutex)
		windows.CloseHandle(mutex)
		runtime.UnlockOSThread()
	}, nil
}
