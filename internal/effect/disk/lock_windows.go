package disk

import (
	"errors"
	"os"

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
