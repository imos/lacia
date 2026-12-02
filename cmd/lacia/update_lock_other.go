//go:build !windows

package main

import (
	"errors"
	"os"

	"github.com/imos/lacia-system/internal/effect/disk"
)

func acquireWindowsInstallLock(*disk.Dir) (*os.File, error) {
	return nil, errors.New("Windowsの試験版のロックはWindowsで使います")
}
