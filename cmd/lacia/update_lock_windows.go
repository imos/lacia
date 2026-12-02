package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/imos/lacia-system/internal/effect/disk"
	"golang.org/x/sys/windows"
)

// Closing the handle releases the lock even after the updater crashes.
func acquireWindowsInstallLock(tools *disk.Dir) (*os.File, error) {
	file, err := tools.OpenLock("install.lock", 0o600)
	if err != nil {
		return nil, err
	}
	var position windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &position); err != nil {
		file.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, errors.New("レイシアの導入または更新が進んでいます。終わってから、もう一度実行してください")
		}
		return nil, fmt.Errorf("導入や更新のためにロックを取れませんでした: %w", err)
	}
	return file, nil
}
