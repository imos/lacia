package platform

import (
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// ExeSuffix ends the file name of a program: Windows runs only the files
// named so, and finds them by the name without it.
const ExeSuffix = ".exe"

// Terminal opens the console of this process, for answers when the
// standard input is something else.
func Terminal() (*os.File, error) { return os.Open("CONIN$") }

// CommandAdvice is the line of PowerShell that puts dir on the PATH of the
// user, for the terminals opened after it.
func CommandAdvice(dir string) string {
	return "[Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';" + dir + "', 'User')"
}

// GuardedFolders are the folders OneDrive syncs: a repository that OneDrive
// and the server both write is known to break, as with iCloud.
func GuardedFolders(string) []Guarded {
	var guarded []Guarded
	seen := map[string]bool{}
	for _, name := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if dir := os.Getenv(name); dir != "" && !seen[dir] {
			seen[dir] = true
			guarded = append(guarded, Guarded{Dir: dir, Why: "OneDriveが同期する場所"})
		}
	}
	return guarded
}

var icu = windows.NewLazySystemDLL("icu.dll")

// TimeZone is the name of the time zone set in Windows, as the records
// keep it (Asia/Tokyo). Windows names zones in its own way (Tokyo Standard
// Time); the ICU that comes with Windows 10 1903 and later translates them.
// It is "" when that cannot be done.
func TimeZone() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\TimeZoneInformation`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	name, _, err := k.GetStringValue("TimeZoneKeyName")
	if err != nil || name == "" || icu.Load() != nil {
		return ""
	}
	convert := icu.NewProc("ucal_getTimeZoneIDForWindowsID")
	if convert.Find() != nil {
		return ""
	}
	key, err := windows.UTF16FromString(name)
	if err != nil {
		return ""
	}
	var id [64]uint16
	var status int32
	// int32_t ucal_getTimeZoneIDForWindowsID(const UChar* winid, int32_t len,
	//     const char* region, UChar* id, int32_t idCapacity, UErrorCode* status)
	length, _, _ := convert.Call(uintptr(unsafe.Pointer(&key[0])), uintptr(len(key)-1), 0,
		uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)), uintptr(unsafe.Pointer(&status)))
	if status > 0 || int32(length) <= 0 || int(int32(length)) > len(id) {
		return ""
	}
	return syscall.UTF16ToString(id[:length])
}
