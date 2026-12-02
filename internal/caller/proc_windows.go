package caller

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func lookup(pid int) (process, error) {
	handle, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return process{}, err
	}
	defer windows.CloseHandle(handle)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(handle, &entry); err == nil; err = windows.Process32Next(handle, &entry) {
		if int(entry.ProcessID) != pid {
			continue
		}
		return process{
			pid: pid, parent: int(entry.ParentProcessID), exe: windows.UTF16ToString(entry.ExeFile[:]),
			started: processStart(entry.ProcessID),
		}, nil
	}
	return process{}, os.ErrNotExist
}

func processStart(pid uint32) int64 {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(handle)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return 0
	}
	return created.Nanoseconds()
}
