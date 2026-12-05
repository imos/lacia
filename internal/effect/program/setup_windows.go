package program

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/sys/windows"
)

func PowerShell() (Program, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return Program{}, fmt.Errorf("Windowsのシステムディレクトリーを取得できませんでした: %w", err)
	}
	return Program{name: filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")}, nil
}

// ShellOpen opens a web page in the default browser. The shell also opens
// files and starts programs by name, so the caller passes only web pages.
func ShellOpen(ctx context.Context, page string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	address, err := windows.UTF16PtrFromString(page)
	if err != nil {
		return err
	}
	open, _ := windows.UTF16PtrFromString("open")
	// Some shell extensions require an STA on the calling thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != syscall.Errno(1) {
		return err
	}
	defer windows.CoUninitialize()
	return windows.ShellExecute(0, open, address, nil, nil, windows.SW_SHOWNORMAL)
}
