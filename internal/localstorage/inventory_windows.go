package localstorage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// openRoot opens each component from its parent, as on Unix, so a link or
// junction on the way is refused rather than followed.
func openRoot(path string) (*os.File, error) {
	volume := filepath.VolumeName(path)
	top := volume + `\`
	handle, err := windows.CreateFile(windows.StringToUTF16Ptr(top), windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: top, Err: err}
	}
	dir := os.NewFile(uintptr(handle), top)
	for name := range strings.SplitSeq(strings.Trim(path[len(volume):], `\`), `\`) {
		if name == "" {
			continue
		}
		next, err := openDir(dir, name)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func openDir(parent *os.File, name string) (*os.File, error) {
	f, err := openAt(parent, name, windows.GENERIC_READ, windows.FILE_DIRECTORY_FILE)
	if err != nil {
		return nil, err
	}
	if stat, err := statOf(f); err != nil || stat.kind != directory {
		f.Close()
		return nil, &os.PathError{Op: "open", Path: f.Name(), Err: errors.New("リンクやジャンクションはたどりません")}
	}
	return f, nil
}

func openFile(parent *os.File, name string) (*os.File, error) {
	return openAt(parent, name, windows.GENERIC_READ, windows.FILE_NON_DIRECTORY_FILE)
}

// openAt opens name in parent's directory itself, not by a path that may
// have changed, and opens a link as itself.
func openAt(parent *os.File, name string, access, options uint32) (*os.File, error) {
	path := filepath.Join(parent.Name(), name)
	object, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	attributes := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(parent.Fd()), ObjectName: object}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, access|windows.SYNCHRONIZE, &attributes, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		options|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_OPEN_FOR_BACKUP_INTENT, 0, 0)
	if ntstatus, ok := err.(windows.NTStatus); ok {
		err = ntstatus.Errno()
	}
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

func statAt(parent *os.File, name string) (node, error) {
	f, err := openAt(parent, name, windows.FILE_READ_ATTRIBUTES, 0)
	if err != nil {
		return node{}, err
	}
	defer f.Close()
	return statOf(f)
}

// fileStandardInfo is FILE_STANDARD_INFO, which x/sys/windows lacks.
type fileStandardInfo struct {
	AllocationSize, EndOfFile int64
	NumberOfLinks             uint32
	DeletePending, Directory  bool
}

func statOf(f *os.File) (node, error) {
	handle := windows.Handle(f.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return node{}, &os.PathError{Op: "stat", Path: f.Name(), Err: err}
	}
	var standard fileStandardInfo
	if err := windows.GetFileInformationByHandleEx(handle, windows.FileStandardInfo, (*byte)(unsafe.Pointer(&standard)), uint32(unsafe.Sizeof(standard))); err != nil {
		return node{}, &os.PathError{Op: "stat", Path: f.Name(), Err: err}
	}
	n := node{
		id:      inode{device: uint64(info.VolumeSerialNumber), number: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)},
		bytes:   standard.AllocationSize,
		updated: time.Unix(0, info.LastWriteTime.Nanoseconds()),
	}
	switch {
	case info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0:
		n.kind = link
	case info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
		n.kind = directory
	}
	return n, nil
}
